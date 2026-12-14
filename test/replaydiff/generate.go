package replaydiff

import (
	"context"
	"hash/fnv"
	"math"
	"math/rand/v2"
	"regexp"
	"regexp/syntax"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/prometheus/prometheus/model/labels"
	"github.com/prometheus/prometheus/promql/parser"
)

// The series a rule is given are made from its selectors and the numbers it
// compares with: a timeline of quiet and active stretches, and for each
// selector a value while quiet and one while active. Choices are tried at
// random (seeded by the rule, so the same every run), each evaluated by
// Prometheus's engine, until the rule's expression returns nothing before
// the first stretch, something through the long one for longer than its
// "for", and nothing again after it.

// tries is how many choices of values are tried for a rule.
const tries = 1500

// maxLookback is the longest a rule may read back for series to be made for
// it, and maxSteps the most evaluations its timeline may take.
const (
	maxLookback = 49 * time.Hour
	maxSteps    = 9000
)

// window is a stretch of the timeline, from the data's start.
type window struct{ from, to time.Duration }

func (w window) in(t time.Duration) bool { return t >= w.from && t < w.to }

// Plan is when a rule's series are active and when the rule is compared.
type Plan struct {
	Every, Sample time.Duration
	// From and End are the period compared, from the data's start.
	From, End time.Duration
	// Active are the stretches the series are active; Dips are moments
	// within them they are quiet again.
	Active, Dips []window
	// Long is the stretch the rule must fire in, and Again where the last
	// one starts.
	Long  window
	Again time.Duration
}

func (p Plan) active(t time.Duration) bool {
	for _, w := range p.Dips {
		if w.in(t) {
			return false
		}
	}
	for _, w := range p.Active {
		if w.in(t) {
			return true
		}
	}
	return false
}

func plan(r Rule, lookback, shortest time.Duration) (Plan, string) {
	e := r.Every()
	if lookback > maxLookback {
		return Plan{}, "it reads more than two days back"
	}
	up := func(d time.Duration) time.Duration { return (d + e - 1) / e * e }
	sample := min(e, 30*time.Second)
	// Four samples at least in the shortest range.
	if shortest > 0 && sample > shortest/4 {
		sample = max(shortest/4, time.Second)
	}
	if lookback >= 6*time.Hour {
		sample = e
	}
	r1, f, k := up(lookback), up(r.For), up(r.Keep)
	p := Plan{Every: e, Sample: sample}
	p.From = up(r1 + f + 10*e + 10*time.Minute)
	at := p.From + 10*e
	short := max(e, up(f/2))
	if f >= 2*e {
		// Too short to fire: its "for" isn't over.
		p.Active = append(p.Active, window{at, at + short})
	}
	at += short + r1 + 5*e
	// Longer than "for" after its dip while pending.
	p.Long = window{at, at + short + f + r1 + 40*e}
	p.Active = append(p.Active, p.Long)
	if f >= 2*e {
		// Quiet once while pending, which starts "for" again.
		p.Dips = append(p.Dips, window{at + short, at + short + e})
	}
	// Quiet twice while firing, for one evaluation and for three.
	p.Dips = append(p.Dips, window{p.Long.to - 20*e, p.Long.to - 19*e}, window{p.Long.to - 12*e, p.Long.to - 9*e})
	p.Again = p.Long.to + r1 + k + 15*e
	p.End = p.Again + f + r1 + 15*e
	p.Active = append(p.Active, window{p.Again, p.End + time.Hour})
	if int(p.End/e) > maxSteps {
		return Plan{}, "its timeline is longer than " + strconv.Itoa(maxSteps) + " evaluations"
	}
	return p, ""
}

// selector is one selector of an expression.
type selector struct {
	name     string
	matchers []*labels.Matcher
	counter  bool
}

func (s selector) key() string {
	m := make([]string, len(s.matchers))
	for i, x := range s.matchers {
		m[i] = x.String()
	}
	slices.Sort(m)
	return strings.Join(m, ",")
}

type analysis struct {
	selectors []selector
	// joined are the labels two sides are matched or grouped by, which every
	// series has.
	joined   []string
	numbers  []float64
	lookback time.Duration
	shortest time.Duration // the shortest range, 0 for none
	clock    bool          // it reads the time
}

func analyze(e parser.Expr) analysis {
	var a analysis
	joined := map[string]bool{"instance": true, "job": true}
	seen := map[string]int{}
	parser.Inspect(e, func(n parser.Node, path []parser.Node) error {
		switch n := n.(type) {
		case *parser.NumberLiteral:
			if !math.IsNaN(n.Val) && !math.IsInf(n.Val, 0) {
				a.numbers = append(a.numbers, n.Val)
			}
		case *parser.StepInvariantExpr:
		case *parser.AggregateExpr:
			if !n.Without {
				for _, l := range n.Grouping {
					joined[l] = true
				}
			}
		case *parser.BinaryExpr:
			if v := n.VectorMatching; v != nil {
				if v.On {
					for _, l := range v.MatchingLabels {
						joined[l] = true
					}
				}
				for _, l := range v.Include {
					joined[l] = true
				}
			}
		case *parser.Call:
			switch n.Func.Name {
			case "time", "timestamp", "hour", "day_of_week", "minute", "month", "year", "day_of_month", "day_of_year", "days_in_month":
				a.clock = true
			case "label_replace", "label_join":
				for i, x := range n.Args {
					if s, ok := x.(*parser.StringLiteral); ok && (n.Func.Name == "label_replace" && i == 3 || n.Func.Name == "label_join" && i >= 3) {
						joined[s.Val] = true
					}
				}
			}
		case *parser.MatrixSelector:
			if a.shortest == 0 || n.Range < a.shortest {
				a.shortest = n.Range
			}
		case *parser.SubqueryExpr:
			if a.shortest == 0 || n.Range < a.shortest {
				a.shortest = n.Range
			}
		case *parser.VectorSelector:
			s := selector{name: n.Name, matchers: n.LabelMatchers}
			back := n.OriginalOffset
			for _, p := range path {
				switch p := p.(type) {
				case *parser.MatrixSelector:
					back += p.Range
				case *parser.SubqueryExpr:
					back += p.Range + p.OriginalOffset
				case *parser.Call:
					switch p.Func.Name {
					case "rate", "irate", "increase", "resets":
						s.counter = true
					}
				}
			}
			a.lookback = max(a.lookback, back)
			if s.name == "" {
				for _, m := range s.matchers {
					if m.Name == labels.MetricName && m.Type == labels.MatchEqual {
						s.name = m.Value
					}
				}
			}
			for _, suffix := range []string{"_total", "_count", "_sum", "_bucket"} {
				s.counter = s.counter || strings.HasSuffix(s.name, suffix)
			}
			if i, ok := seen[s.key()]; ok {
				a.selectors[i].counter = a.selectors[i].counter || s.counter
				return nil
			}
			seen[s.key()] = len(a.selectors)
			a.selectors = append(a.selectors, s)
		}
		return nil
	})
	delete(joined, labels.MetricName)
	delete(joined, "le")
	for l := range joined {
		a.joined = append(a.joined, l)
	}
	slices.Sort(a.joined)
	return a
}

// example is a string a regular expression matches, "" when none is found.
func example(re *syntax.Regexp) string {
	switch re.Op {
	case syntax.OpLiteral:
		return string(re.Rune)
	case syntax.OpCharClass:
		if len(re.Rune) > 0 {
			for i := 0; i+1 < len(re.Rune); i += 2 {
				for _, c := range []rune{'a', 'x', '1', '5', '0'} {
					if c >= re.Rune[i] && c <= re.Rune[i+1] {
						return string(c)
					}
				}
			}
			return string(re.Rune[0])
		}
	case syntax.OpAnyChar, syntax.OpAnyCharNotNL:
		return "0"
	case syntax.OpCapture, syntax.OpPlus:
		return example(re.Sub[0])
	case syntax.OpRepeat:
		return strings.Repeat(example(re.Sub[0]), re.Min)
	case syntax.OpConcat:
		var b strings.Builder
		for _, s := range re.Sub {
			b.WriteString(example(s))
		}
		return b.String()
	case syntax.OpAlternate:
		return example(re.Sub[0])
	}
	return ""
}

// valueFor is a value the matchers of one label all match, def when it does.
func valueFor(ms []*labels.Matcher, def string) (string, bool) {
	candidates := []string{def}
	for _, m := range ms {
		switch m.Type {
		case labels.MatchEqual:
			candidates = append(candidates, m.Value)
		case labels.MatchRegexp:
			if re, err := syntax.Parse(m.Value, syntax.Perl); err == nil {
				candidates = append(candidates, example(re))
				if re.Op == syntax.OpAlternate {
					for _, s := range re.Sub {
						candidates = append(candidates, example(s))
					}
				}
			}
			candidates = append(candidates, strings.Split(regexp.MustCompile(`[()^$]`).ReplaceAllString(m.Value, ""), "|")...)
		}
	}
	candidates = append(candidates, "other", "1", "0", "200", "true", "")
next:
	for _, c := range candidates {
		for _, m := range ms {
			if !m.Matches(c) {
				continue next
			}
		}
		return c, true
	}
	return "", false
}

// entities name the sets of series a selector gets, each a little after the
// one before.
var entities = []string{"a", "b", "c", "d", "e"}

// variant is how a try's entities are told apart.
type variant struct {
	// n is how many entities there are; still has all but the first stay
	// quiet.
	n     int
	still bool
	// same are the labels every entity has one value of; instance never is.
	same map[string]bool
	// shared has every selector carry the labels another's matchers pin, as
	// the metrics of one exporter do.
	shared bool
}

// variant is the try-th choice: two entities told apart by every label
// first, then at random.
func (a analysis) variant(r *rand.Rand, try int) variant {
	v := variant{n: 2, same: map[string]bool{}, shared: try%2 == 1}
	if try < 2*len(fixed) {
		return v
	}
	v.n = pick(r, []int{2, 2, 2, 3, 3, 5})
	v.still = r.IntN(4) == 0
	v.shared = r.IntN(2) == 0
	all := r.IntN(3)
	for _, l := range a.joined {
		v.same[l] = l != "instance" && (all == 1 || all == 2 && r.IntN(2) == 0)
	}
	return v
}

// seriesLabels are the label sets of one selector for one entity: one, or
// one a bucket of a histogram.
func (a analysis) seriesLabels(s selector, entity string, v variant) ([]labels.Labels, bool) {
	by := map[string][]*labels.Matcher{}
	for _, m := range s.matchers {
		by[m.Name] = append(by[m.Name], m)
	}
	// What other selectors pin a joined label to, so that the sides match.
	pinned := map[string]string{}
	for _, o := range a.selectors {
		for _, m := range o.matchers {
			if m.Name != labels.MetricName && (m.Type == labels.MatchEqual || m.Type == labels.MatchRegexp) {
				if v, ok := valueFor([]*labels.Matcher{m}, ""); ok && v != "" {
					if _, has := pinned[m.Name]; !has {
						pinned[m.Name] = v
					}
				}
			}
		}
	}
	name := s.name
	if name == "" {
		v, ok := valueFor(by[labels.MetricName], "made_up_metric")
		if !ok {
			return nil, false
		}
		name = v
	}
	m := map[string]string{labels.MetricName: name}
	suffix := func(l string) string {
		if v.same[l] {
			return entities[0]
		}
		return entity
	}
	for _, l := range a.joined {
		def := l + "-" + suffix(l)
		if p, ok := pinned[l]; ok && l != "instance" {
			def = p
		}
		m[l] = def
	}
	if v.shared {
		for _, o := range a.selectors {
			for _, x := range o.matchers {
				if x.Name == labels.MetricName || x.Name == "le" || x.Name == "instance" {
					continue
				}
				if _, has := m[x.Name]; !has {
					m[x.Name] = x.Name + "-" + suffix(x.Name)
				}
			}
		}
		for l, p := range pinned {
			if l != "le" && l != "instance" {
				m[l] = p
			}
		}
	}
	for l, ms := range by {
		if l == labels.MetricName || l == "le" {
			continue
		}
		def := l + "-" + suffix(l)
		if have, ok := m[l]; ok {
			def = have
		}
		value, ok := valueFor(ms, def)
		if !ok {
			return nil, false
		}
		m[l] = value
	}
	les := []string{}
	if ms := by["le"]; ms != nil {
		le, ok := valueFor(ms, "+Inf")
		if !ok {
			return nil, false
		}
		m["le"] = le
	} else if strings.HasSuffix(name, "_bucket") {
		les = a.buckets()
	}
	if len(les) == 0 {
		return []labels.Labels{labels.FromMap(m)}, true
	}
	var out []labels.Labels
	for _, le := range les {
		m["le"] = le
		out = append(out, labels.FromMap(m))
	}
	return out, true
}

// buckets are a histogram's bounds: the usual ones, and past each number the
// expression compares with, so that a quantile can come to more than it.
func (a analysis) buckets() []string {
	bounds := []float64{0.005, 0.05, 0.25, 1, 5, 30}
	for _, n := range a.numbers {
		if n > 0 {
			bounds = append(bounds, n, n*4)
		}
	}
	slices.Sort(bounds)
	var out []string
	for _, b := range slices.Compact(bounds) {
		out = append(out, strconv.FormatFloat(b, 'g', -1, 64))
	}
	return append(out, "+Inf")
}

// The kinds of value a selector's series take.
const (
	gauge    = iota // a level while quiet and one while active
	counter         // a rate while quiet and one while active, summed from base
	clock           // the time, and what is added to it while quiet and active
	flapping        // gauge, the two levels by turns while active
)

type shape struct {
	kind                  int
	base, quiet, active   float64
	noneQuiet, noneActive bool
	// bucket is the first bucket of a histogram that counts.
	bucket int
}

func (s shape) values(p Plan, start time.Time, offset time.Duration, bucket int) ([]float64, []bool) {
	n := int((p.End+p.Every)/p.Sample) + 1
	vs, gone := make([]float64, n), make([]bool, n)
	sum := s.base
	for i := range n {
		t := time.Duration(i) * p.Sample
		on := p.active(t - offset)
		v, none := s.quiet, s.noneQuiet
		if on {
			v, none = s.active, s.noneActive
		}
		switch s.kind {
		case counter:
			if bucket >= 0 && bucket < s.bucket {
				v = 0
			}
			sum += v * p.Sample.Seconds()
			v = sum
		case clock:
			v += float64(start.Add(t).Unix())
		case flapping:
			if on && i%2 == 1 {
				v = s.quiet
			}
		}
		vs[i], gone[i] = v, none
	}
	return vs, gone
}

func (a analysis) levels() []float64 {
	out := []float64{0, 1, 1, 0, 2, -1, 5, 10, 50, 100, 1000, 1e6, 1e9, 1e12}
	for _, n := range a.numbers {
		out = append(out, n, n*0.5, n*2, n+1, n-1, n*1.01, n*0.99, 1-n)
	}
	return out
}

func (a analysis) rates() []float64 {
	out := []float64{0, 0, 0.001, 0.01, 0.1, 1, 1, 10, 100, 1000, 1e6, 1e9}
	for _, n := range a.numbers {
		if n > 0 {
			out = append(out, n, n*2, n/2)
		}
	}
	return out
}

func pick[T any](r *rand.Rand, of []T) T { return of[r.IntN(len(of))] }

// fixed are the levels or rates tried first, for every selector alike.
var fixed = []struct{ q, a float64 }{{0, 1}, {1, 0}, {0, 100}, {100, 0}, {0, 1e12}, {1, 1}}

// shapes is the try-th choice of a shape for each selector.
func (a analysis) shapes(r *rand.Rand, try int) []shape {
	levels, rates := a.levels(), a.rates()
	offsets := []float64{-1e8, -40 * 86400, -86400, -7200, -600, -60, 0, 60, 600, 7200, 86400, 1e8}
	for _, n := range a.numbers {
		offsets = append(offsets, n*2, -n*2, n/2, -n/2)
		// Seconds compared in hours or days.
		for _, unit := range []float64{3600, 86400} {
			if math.Abs(n) < 1000 {
				offsets = append(offsets, (n+1)*unit, (n-1)*unit, -(n+1)*unit)
			}
		}
	}
	out := make([]shape, len(a.selectors))
	for i, s := range a.selectors {
		sh := shape{kind: gauge, bucket: r.IntN(len(a.buckets()))}
		if s.counter {
			sh.kind = counter
		}
		switch {
		case try < 2*len(fixed):
			sh.quiet, sh.active = fixed[try/2].q, fixed[try/2].a
			sh.bucket = len(a.buckets()) - 1
		default:
			switch x := r.IntN(100); {
			case a.clock && x < 40:
				sh.kind = clock
			case x < 48:
				sh.kind = flapping
			case x < 58:
				sh.kind = gauge
			case x < 68:
				sh.kind = counter
			}
			switch sh.kind {
			case counter:
				sh.quiet, sh.active = pick(r, rates), pick(r, rates)
				sh.base = pick(r, []float64{0, 0, 0, 100, 1e6, 1e9, 1e12})
				if sh.base > 0 && r.IntN(3) == 0 {
					sh.active = -sh.active
				}
			case clock:
				sh.quiet, sh.active = pick(r, offsets), pick(r, offsets)
			default:
				sh.quiet, sh.active = pick(r, levels), pick(r, levels)
			}
			switch r.IntN(20) {
			case 0:
				sh.noneQuiet = true
			case 1:
				sh.noneActive = true
			}
		}
		out[i] = sh
	}
	return out
}

// Generated are the series made for a rule.
type Generated struct {
	Data *Data
	Plan Plan
	// Resolves says the expression returned nothing again after the long
	// stretch; a rule that only ever begins to hold has false.
	Resolves bool
}

// Generate makes series a rule fires and resolves over, or says why it
// couldn't.
func Generate(ctx context.Context, r Rule) (*Generated, string) {
	expr, err := promParser.ParseExpr(r.Expr)
	if err != nil {
		return nil, "Prometheus's parser refuses it: " + err.Error()
	}
	a := analyze(expr)
	p, why := plan(r, a.lookback, a.shortest)
	if why != "" {
		return nil, why
	}
	// A moment of a Wednesday at noon, on the evaluations' own grid.
	start := time.Date(2026, 3, 4, 12, 0, 0, 0, time.UTC).Truncate(p.Every)
	h := fnv.New64a()
	h.Write([]byte(r.Expr))
	rnd := rand.New(rand.NewPCG(h.Sum64(), 1))
	engine := engine(p.Every)
	n := tries
	if len(a.selectors) == 0 {
		n = 1
	}
	var partial *Generated
	for try := range n {
		v := a.variant(rnd, try)
		shapes := a.shapes(rnd, try)
		d := &Data{Start: start, Every: p.Sample}
		seen := map[uint64]bool{}
		for i, sel := range a.selectors {
			for e := range v.n {
				ls, ok := a.seriesLabels(sel, entities[e], v)
				if !ok {
					return nil, "no labels match its selector {" + sel.key() + "}"
				}
				for _, l := range ls {
					if seen[l.Hash()] {
						continue
					}
					seen[l.Hash()] = true
					b := -1
					if le := l.Get("le"); le != "" {
						b = slices.Index(a.buckets(), le)
					}
					offset := time.Duration(e) * 3 * p.Every
					if v.still && e > 0 {
						offset = 100 * 24 * time.Hour // never active
					}
					vs, gone := shapes[i].values(p, start, offset, b)
					d.Series = append(d.Series, Series{Labels: l, Values: vs, Missing: gone})
				}
			}
		}
		m, err := d.Range(ctx, engine, r.Expr, start, start.Add(p.End), p.Every)
		if err != nil {
			continue
		}
		if len(a.selectors) == 0 {
			if len(m) > 0 {
				return &Generated{Data: d, Plan: p}, ""
			}
			break
		}
		// Held by one label set for long enough to fire: what only one or
		// another holds at each moment never does.
		early, ran, resolves := false, false, false
		need := int((r.For+p.Every-1)/p.Every) + 3
		for _, s := range m {
			held := make([]bool, int(p.End/p.Every)+1)
			for _, pt := range s.Floats {
				held[int((pt.T-start.UnixMilli())/p.Every.Milliseconds())] = true
			}
			early = early || slices.Contains(held[:int(p.From/p.Every)+5], true)
			run, fired := 0, false
			for i := int(p.Long.from / p.Every); i < int(p.Again/p.Every); i++ {
				if held[i] {
					run++
					fired = fired || run >= need
				} else {
					run = 0
					resolves = resolves || fired
				}
			}
			ran = ran || fired
		}
		if early {
			continue
		}
		switch {
		case ran && resolves:
			return &Generated{Data: d, Plan: p, Resolves: true}, ""
		case ran && partial == nil:
			partial = &Generated{Data: d, Plan: p}
		}
	}
	if partial != nil {
		return partial, ""
	}
	return nil, "no values tried make it fire"
}
