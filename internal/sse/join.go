package sse

import (
	"context"
	bin "encoding/binary"
	"errors"
	"fmt"
	"hash/maphash"
	"maps"
	"slices"
	"strconv"
	"strings"
)

// DefaultItems is the most items one evaluation's math may make, steps
// together, unless Limits says otherwise: a tenth of --max-samples at its
// default.
const DefaultItems = 1_000_000

// MinItems is the least the bound is ever set to, whatever --max-samples
// is.
const MinItems = 100_000

// ItemsFor is the bound on one evaluation's math for a --max-samples: a
// tenth of it, never fewer than MinItems.
func ItemsFor(maxSamples int) int { return max(maxSamples/10, MinItems) }

// DefaultGrafanaBytes is Grafana's own limit on a math step's memory
// ([expressions] math_expression_memory_limit): 1 GiB.
const DefaultGrafanaBytes int64 = 1 << 30

// Limits are what the math of one evaluation may cost.
type Limits struct {
	// Items is Lapilli's own bound: the most items the steps of one
	// evaluation's math make together, the pairs they give, and the
	// lookups and group comparisons it takes to find them. 0 is
	// DefaultItems.
	Items int
	// GrafanaBytes is Grafana's limit on a step's estimated memory
	// (--grafana-math-limit); 0 for none.
	GrafanaBytes int64
	// Points says, of a ref the math reads, how many points each of its
	// series has in Grafana when it is an unreduced range query (series, to
	// Grafana's math), and 0 when it is a number. nil is 0 for every ref.
	Points func(ref string) int
	// Ctx, when set, is looked at as the math's work is charged (every
	// checkEvery units), so that a backtest that has timed out stops in the
	// middle of a heavy evaluation, not after it. The error is Ctx.Err().
	Ctx context.Context
}

// checkEvery is how many units of charge pass between two looks at the
// context.
const checkEvery = 4096

// bytesPerUnit is how many bytes of labels a join hashes or compares for
// one unit of charge, beyond the first bytesPerUnit of each, which the
// series' own unit pays: a label set under two of them costs nothing more,
// so an ordinary rule is charged as it always was.
const bytesPerUnit = 1024

// A Run is one evaluation's math: the steps of one or more expressions
// worked out at one evaluation time, which together keep to its Limits.
type Run struct {
	lim  Limits
	seed maphash.Seed
	used int
	cur  Expr // the step being joined, for the errors
	// walked is how many entries of an index's buckets the joins have
	// looked at (each charged to used before it is, but for the first of
	// each, which its lane's unit pays).
	walked int
	// next is the charge at which the context is looked at next.
	next int
	// ptsL and ptsR are the points of a series on each side of the step
	// being joined, in Grafana's estimate of it; 0 for a side of numbers.
	ptsL, ptsR int
}

// NewRun starts the math of an evaluation.
func NewRun(l Limits) *Run {
	if l.Items <= 0 {
		l.Items = DefaultItems
	}
	return &Run{lim: l}
}

// ErrTooMany is what a step gives when the math of one evaluation is past
// Lapilli's own bound: errors.Is finds it in a *TooManyError.
var ErrTooMany = errors.New("the math of one evaluation is more than Lapilli works out")

// TooManyError says which step of the math went past the bound, and how
// many series each of its sides had.
type TooManyError struct {
	Step        string
	Left, Right int
	Bound       int
}

func (e *TooManyError) Error() string {
	return fmt.Sprintf("%s: more than %d items (a tenth of --max-samples, at least %d) at the step %s, with %d series on its left and %d on its right",
		ErrTooMany.Error(), e.Bound, MinItems, e.Step, e.Left, e.Right)
}

func (e *TooManyError) Unwrap() error { return ErrTooMany }

// A GrafanaError is an evaluation Grafana itself ends in an Error: the
// replay does what the rule's execErrState says at it.
type GrafanaError interface {
	error
	grafanaError()
}

// IsGrafanaError reports whether err is one Grafana would have too.
func IsGrafanaError(err error) bool {
	var g GrafanaError
	return errors.As(err, &g)
}

// LimitError is a step past Grafana's memory limit.
type LimitError struct {
	Step  string
	Limit int64
}

func (e *LimitError) Error() string {
	return fmt.Sprintf("its math step %s is estimated at more than the %d bytes of Grafana's math limit (--grafana-math-limit)", e.Step, e.Limit)
}
func (*LimitError) grafanaError() {}

// RepeatedError is a condition that gives two results of the same labels.
type RepeatedError struct{ Labels map[string]string }

func (e *RepeatedError) Error() string {
	return "its condition gives two results labelled " + FormatLabels(e.Labels)
}
func (*RepeatedError) grafanaError() {}

// FormatLabels writes a label set as {pod="a", ns="b"}, names in order.
func FormatLabels(l map[string]string) string {
	var b strings.Builder
	b.WriteByte('{')
	for i, k := range slices.Sorted(maps.Keys(l)) {
		if i > 0 {
			b.WriteString(", ")
		}
		b.WriteString(k + "=" + strconv.Quote(l[k]))
	}
	b.WriteByte('}')
	return b.String()
}

// Repeated finds, in the results of a condition, two of the same labels,
// which Grafana can't tell apart and ends the evaluation in an Error on.
func Repeated(s Set) (map[string]string, bool) {
	seen := make(map[string]struct{}, len(s))
	for _, it := range s {
		k := it.key()
		if _, dup := seen[k]; dup {
			return it.Labels, true
		}
		seen[k] = struct{}{}
	}
	return nil, false
}

// Per pair, Grafana estimates a step's memory as the labels' bytes and
// this much besides; with series on a side, also pointBytes a point, and
// bothSeriesBytes more when both sides are series (states.md, section 6).
const (
	pairBytes       = 500
	pointBytes      = 40
	bothSeriesBytes = 88
)

// Points is how many points a series of e's result has in Grafana, as the
// refs it reads do (of): the most of its inputs', 0 for numbers.
func Points(e Expr, of func(ref string) int) int {
	if of == nil {
		return 0
	}
	switch e := e.(type) {
	case ref:
		return of(string(e))
	case unaryOp:
		return Points(e.e, of)
	case call:
		return Points(e.arg, of)
	case binary:
		return max(Points(e.l, of), Points(e.r, of))
	}
	return 0
}

// group is the items of a side with the same names of labels, by index.
type group struct {
	names []string
	items []int
}

func namesKey(names []string) string { return keyOf(names, nil) }

// groupsOf sorts a side's items by their names of labels, in the order
// each set of names first appears.
func groupsOf(s Set) []*group {
	var out []*group
	by := map[string]*group{}
	for i, it := range s {
		names := slices.Sorted(maps.Keys(it.Labels))
		k := namesKey(names)
		g := by[k]
		if g == nil {
			g = &group{names: names}
			by[k] = g
			out = append(out, g)
		}
		g.items = append(g.items, i)
	}
	return out
}

// Relations of one group's names to another's.
const (
	apart = iota // neither has the other's: their series never pair
	equal
	moreNames // the left's names include the right's, and more
	fewerNames
)

func relation(a, b []string) int {
	switch {
	case slices.Equal(a, b):
		return equal
	case len(a) > len(b) && within(b, a):
		return moreNames
	case len(a) < len(b) && within(a, b):
		return fewerNames
	}
	return apart
}

// within reports whether every name of small (sorted) is in big (sorted).
func within(small, big []string) bool {
	i := 0
	for _, n := range big {
		if i < len(small) && small[i] == n {
			i++
		}
	}
	return i == len(small)
}

// sameCut reports whether two label sets agree on every one of names.
func sameCut(a, b map[string]string, names []string) bool {
	for _, k := range names {
		if a[k] != b[k] {
			return false
		}
	}
	return true
}

func labelBytes(l map[string]string) int64 {
	n := int64(0)
	for k, v := range l {
		n += int64(len(k) + len(v))
	}
	return n
}

// pairing is one pair of the join: the left item, the right, and whether
// the pair takes the right's labels (it has more of them).
type pairing struct {
	l, r  int32
	right bool
}

// stepText is the step being joined, as written, cut to 80 bytes.
func (r *Run) stepText() string {
	if r.cur == nil {
		return ""
	}
	step := Format(r.cur)
	if len(step) > 80 {
		step = step[:77] + "..."
	}
	return step
}

func (r *Run) tooMany(nl, nr int) error {
	return &TooManyError{Step: r.stepText(), Left: nl, Right: nr, Bound: r.lim.Items}
}

// charge counts n more items, lookups or comparisons of the evaluation's
// math, and fails once it is past its bound.
func (r *Run) charge(n, nl, nr int) error {
	r.used += n
	if r.used > r.lim.Items {
		return r.tooMany(nl, nr)
	}
	if r.lim.Ctx != nil && r.used >= r.next {
		r.next = r.used + checkEvery
		return r.lim.Ctx.Err()
	}
	return nil
}

// cutBytes is the bytes of the names and values of lbl that a cut to names
// holds: what hashing or comparing it reads.
func cutBytes(lbl map[string]string, names []string) int {
	n := 0
	for _, k := range names {
		n += len(k) + len(lbl[k])
	}
	return n
}

// chargeBytes counts what reading n bytes of labels costs beyond the unit
// of the series that holds them: one unit for each whole bytesPerUnit past
// the first.
func (r *Run) chargeBytes(n, nl, nr int) error {
	if u := n/bytesPerUnit - 1; u > 0 {
		return r.charge(u, nl, nr)
	}
	return nil
}

// Charge counts the n items a step makes without pairing (a function, a
// negation, a threshold, a reduce, a comparison made to say 1 or 0) against
// the run's bound, before it makes them, so that a chain of such steps is
// refused at the bound as a chain of joins is. step is the step as it is
// written, for the error; in is how many series it reads.
func (r *Run) Charge(n int, step string, in int) error {
	r.used += n
	if r.used > r.lim.Items {
		if len(step) > 80 {
			step = step[:77] + "..."
		}
		return &TooManyError{Step: step, Left: in, Bound: r.lim.Items}
	}
	return nil
}

// chargeStep is Charge for the expression being worked out.
func (r *Run) chargeStep(e Expr, in int) error {
	if r == nil {
		return nil
	}
	r.cur = e
	return r.Charge(in, r.stepText(), in)
}

// Join pairs two sets as Grafana's math does, with the limits of no run
// in particular (Limits{}): see Run.Join.
func Join(l, r Set, f func(x, y float64) float64) (Set, error) {
	return NewRun(Limits{}).Join(l, r, f)
}

// Join pairs two sets the way Grafana's math does:
//
//   - a side with nothing gives nothing;
//   - each series of the left meets each of the right, in that order, and
//     they pair when their labels are equal, or either has none (the pair
//     takes the other's), or one's contain the other's (the pair takes the
//     bigger's); two of as many labels that differ never pair;
//   - when nothing paired and each side is one series, the two pair anyway,
//     with no labels;
//   - repeats are kept.
//
// The pairs are found by index, not by meeting each with each: the series of
// a side are grouped by their names of labels, and a group can pair only
// with one whose names are the same, fewer or more. The work is counted,
// with the pairs it makes, against the run's bound (Limits.Items); and,
// before any pair is made, a step's memory is estimated as Grafana
// estimates it, and past Grafana's limit the step is its Error.
func (r *Run) Join(l, rt Set, f func(x, y float64) float64) (Set, error) {
	if len(l) == 0 || len(rt) == 0 {
		return nil, nil
	}
	nl, nr := len(l), len(rt)
	if err := r.charge(nl+nr, nl, nr); err != nil {
		return nil, err
	}
	gl, gr := groupsOf(l), groupsOf(rt)
	// For each group of the left, the groups of the right it can pair
	// with, and how to find its partners in each. Lanes that cut a right
	// group to the same names share one index of it, and an index holds the
	// positions of the right's items under a 64-bit hash of their labels cut
	// to those names (a hit is checked against the labels), so what a lane
	// costs in memory is what it was charged, not the size of the labels.
	type index struct {
		names  []string
		byHash map[uint64][]int
	}
	type lane struct {
		g    *group
		rel  int
		idx  *index
		slot int // which of the left group's cuts is this lane's
	}
	type cutKeyOf struct {
		g    int
		cuts string
	}
	indexes := map[cutKeyOf]*index{}
	var h maphash.Hash
	if r.seed == (maphash.Seed{}) {
		r.seed = maphash.MakeSeed()
	}
	h.SetSeed(r.seed)
	// Each name and value is written after its length, so that no label
	// set's bytes are another's whatever its values hold: sets made to
	// share a hash would otherwise share a bucket.
	var lenBuf [bin.MaxVarintLen64]byte
	writeLen := func(n int) { h.Write(lenBuf[:bin.PutUvarint(lenBuf[:], uint64(n))]) }
	hashCut := func(lbl map[string]string, names []string) (uint64, error) {
		// What is hashed is charged before it is: a label of a megabyte
		// costs a thousand units a time it is hashed.
		if err := r.chargeBytes(cutBytes(lbl, names), nl, nr); err != nil {
			return 0, err
		}
		h.Reset()
		for _, k := range names {
			writeLen(len(k))
			h.WriteString(k)
			v := lbl[k]
			writeLen(len(v))
			h.WriteString(v)
		}
		return h.Sum64(), nil
	}
	lanes := make([][]lane, len(gl))
	cutsOf := make([][][]string, len(gl)) // per left group, the distinct cut names of its lanes
	for i, a := range gl {
		slots := map[string]int{}
		for bi, b := range gr {
			if err := r.charge(1+len(a.names)+len(b.names), nl, nr); err != nil {
				return nil, err
			}
			rel := relation(a.names, b.names)
			if rel == apart {
				continue
			}
			cut := a.names
			if rel == moreNames {
				cut = b.names
			}
			ck := namesKey(cut)
			slot, ok := slots[ck]
			if !ok {
				slot = len(cutsOf[i])
				slots[ck] = slot
				cutsOf[i] = append(cutsOf[i], cut)
			}
			ix := indexes[cutKeyOf{bi, ck}]
			if ix == nil {
				// The right's items are keyed by their labels cut to the
				// names of the side with fewer.
				if err := r.charge(len(b.items), nl, nr); err != nil {
					return nil, err
				}
				ix = &index{names: cut, byHash: make(map[uint64][]int, len(b.items))}
				for _, j := range b.items {
					hv, err := hashCut(rt[j].Labels, cut)
					if err != nil {
						return nil, err
					}
					ix.byHash[hv] = append(ix.byHash[hv], j)
				}
				indexes[cutKeyOf{bi, ck}] = ix
			}
			lanes[i] = append(lanes[i], lane{g: b, rel: rel, idx: ix, slot: slot})
		}
	}
	groupOf := make([]int, len(l))
	for i, g := range gl {
		for _, it := range g.items {
			groupOf[it] = i
		}
	}
	var pairs []pairing
	var est int64
	var hs []uint64
	var cb []int // the bytes of each of the left item's cuts
	for i := range l {
		ls := lanes[groupOf[i]]
		cuts := cutsOf[groupOf[i]]
		// Every lane walked is work, and counted (a cut hashed is one of them:
		// there are no more cuts than lanes).
		if err := r.charge(1+len(ls), nl, nr); err != nil {
			return nil, err
		}
		a := l[i]
		hs, cb = hs[:0], cb[:0]
		for _, c := range cuts {
			hv, err := hashCut(a.Labels, c)
			if err != nil {
				return nil, err
			}
			hs = append(hs, hv)
			cb = append(cb, cutBytes(a.Labels, c))
		}
		var cand []int
		var from []int
		for n, ln := range ls {
			var js []int
			// Walking a bucket is work, counted before it is done: the
			// first entry is what the lane's own unit pays (a well-formed
			// pairing has one), each more is a unit; and each entry
			// compared is the cut's bytes read again.
			bucket := ln.idx.byHash[hs[ln.slot]]
			if len(bucket) > 0 {
				if err := r.charge(len(bucket)-1, nl, nr); err != nil {
					return nil, err
				}
				if extra := cb[ln.slot]/bytesPerUnit - 1; extra > 0 {
					if err := r.charge(len(bucket)*extra, nl, nr); err != nil {
						return nil, err
					}
				}
			}
			r.walked += len(bucket)
			for _, j := range bucket {
				if sameCut(a.Labels, rt[j].Labels, ln.idx.names) {
					js = append(js, j)
				}
			}
			if len(ls) == 1 {
				cand = js
				break
			}
			cand = append(cand, js...)
			for range js {
				from = append(from, n)
			}
		}
		if len(ls) > 1 {
			order := make([]int, len(cand))
			for n := range order {
				order[n] = n
			}
			slices.SortFunc(order, func(x, y int) int { return cand[x] - cand[y] })
			sorted := make([]int, len(cand))
			rels := make([]int, len(cand))
			for n, o := range order {
				sorted[n], rels[n] = cand[o], ls[from[o]].rel
			}
			cand = sorted
			for n, j := range cand {
				var err error
				if pairs, est, err = r.pair(pairs, est, l, rt, i, j, rels[n] == fewerNames); err != nil {
					return nil, err
				}
			}
			continue
		}
		for _, j := range cand {
			var err error
			if pairs, est, err = r.pair(pairs, est, l, rt, i, j, ls[0].rel == fewerNames); err != nil {
				return nil, err
			}
		}
	}
	if len(pairs) == 0 && nl == 1 && nr == 1 {
		a, b := l[0], rt[0]
		if a.Pts == nil && b.Pts == nil {
			return Set{{V: f(a.V, b.V)}}, nil
		}
		// The pair Grafana makes of one series a side that matched
		// nothing is estimated like any other (estimateBinaryMemory).
		if _, err := r.estimate(0, a, b, nil); err != nil {
			return nil, err
		}
		pts, err := r.pairPoints(a, b, f, nl, nr)
		if err != nil {
			return nil, err
		}
		return Set{{Pts: pts}}, nil
	}
	out := make(Set, len(pairs))
	for n, p := range pairs {
		a, b := l[p.l], rt[p.r]
		it := Item{Labels: a.Labels, Key: a.Key}
		if p.right {
			it = Item{Labels: b.Labels, Key: b.Key}
		}
		if a.Pts == nil && b.Pts == nil {
			it.V = f(a.V, b.V)
		} else {
			var err error
			if it.Pts, err = r.pairPoints(a, b, f, nl, nr); err != nil {
				return nil, err
			}
		}
		out[n] = it
	}
	return out, nil
}

// pair adds the pair of left item i and right item j, counting it against
// the bound and, with its estimated memory, against Grafana's limit.
func (r *Run) pair(pairs []pairing, est int64, l, rt Set, i, j int, right bool) ([]pairing, int64, error) {
	pick := l[i]
	if right {
		pick = rt[j]
	}
	est, err := r.estimate(est, l[i], rt[j], pick.Labels)
	if err != nil {
		return nil, 0, err
	}
	if err := r.charge(1, len(l), len(rt)); err != nil {
		return nil, 0, err
	}
	return append(pairs, pairing{int32(i), int32(j), right}), est, nil
}

// estimate adds the memory Grafana estimates for the pair a, b to est
// (estimateBinaryMemory, pkg/expr/mathexp/exp.go, v13.3.2) and fails past
// its limit: the labels' bytes (of the pair's, labels, for items that are
// numbers) and 500, and for the output series, as long as the longer of the
// two, 40 bytes a point and 88 a point more when both have points. The points are those the items carry; items that carry none are a
// side the refs' points say (Limits.Points), 40 bytes a point of the longest
// and 88 a point more when both sides have some (pairCost's outputDP times
// bytesPerBPoint).
func (r *Run) estimate(est int64, a, b Item, labels map[string]string) (int64, error) {
	if a.Pts == nil && b.Pts == nil {
		est += labelBytes(labels) + pairBytes
		if pts := int64(max(r.ptsL, r.ptsR)); pts > 0 {
			est += pointBytes * pts
			if r.ptsL > 0 && r.ptsR > 0 {
				est += bothSeriesBytes * pts
			}
		}
	} else {
		na, nb := int64(a.Pts.Len()), int64(b.Pts.Len())
		out := max(na, nb)
		est += max(labelBytes(a.Labels), labelBytes(b.Labels)) + pairBytes + out*pointBytes
		if na > 0 && nb > 0 {
			est += out * bothSeriesBytes
		}
	}
	if r.lim.GrafanaBytes > 0 && est > r.lim.GrafanaBytes {
		return 0, &LimitError{Step: r.stepText(), Limit: r.lim.GrafanaBytes}
	}
	return est, nil
}
