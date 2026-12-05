package sse

// Samples is a series' points through time, as Grafana's math sees a range
// query: times in milliseconds (a time is the same time to the math when it
// is the same millisecond, as both data sources' answers are read to it) and
// a value for each, in the order the series has them.
//
// An Item holds a *Samples rather than the slices, or a value of it: the math
// of an evaluation makes items in the millions, nearly all of them numbers,
// and a pointer is 8 bytes where two slices would be 48 on each.
type Samples struct {
	T []int64
	V []float64
}

// Len is how many points p has; a nil p has none.
func (p *Samples) Len() int {
	if p == nil {
		return 0
	}
	return len(p.T)
}

// mapPoints works f out at each point of p, the times kept (Grafana's
// unarySeries, and a function over a series). A look at each point and each
// point made are charged before they are done; n is how many series the step
// has, for its error.
func (r *Run) mapPoints(p *Samples, f func(float64) float64, n int) (*Samples, error) {
	if err := r.charge(2*len(p.T), n, 0); err != nil {
		return nil, err
	}
	out := &Samples{T: append([]int64(nil), p.T...), V: make([]float64, len(p.V))}
	for i, v := range p.V {
		out.V[i] = f(v)
	}
	return out, nil
}

// Map works f out at each point of p, the times kept, as a threshold's
// predicate or a function is over a series: each point looked at and made is
// charged to the run before it is done. n is how many series the step has,
// for the error.
func (r *Run) Map(p *Samples, f func(float64) float64, n int) (*Samples, error) {
	return r.mapPoints(p, f, n)
}

// seriesNumber works f out at each point of s with a number, which is f's
// left argument when numberFirst (Grafana's biSeriesNumber), the times kept.
func (r *Run) seriesNumber(s *Samples, v float64, numberFirst bool, f func(x, y float64) float64, nl, nr int) (*Samples, error) {
	if err := r.charge(2*len(s.T), nl, nr); err != nil {
		return nil, err
	}
	out := &Samples{T: append([]int64(nil), s.T...), V: make([]float64, len(s.V))}
	for i, x := range s.V {
		if numberFirst {
			out.V[i] = f(v, x)
		} else {
			out.V[i] = f(x, v)
		}
	}
	return out, nil
}

// seriesSeries pairs two series by time as Grafana's biSeriesSeries does:
// the points whose time both have, in a's order and at a's times; a time
// either lacks is dropped, and of a time b has twice the last is the one
// found (Grafana keeps b's points in a map). Each point of b indexed, each
// of a looked up, and each point made is charged before it is done.
func (r *Run) seriesSeries(a, b *Samples, f func(x, y float64) float64, nl, nr int) (*Samples, error) {
	if err := r.charge(len(a.T)+len(b.T), nl, nr); err != nil {
		return nil, err
	}
	at := make(map[int64]float64, len(b.T))
	for i, t := range b.T {
		at[t] = b.V[i]
	}
	out := &Samples{}
	for i, t := range a.T {
		bv, ok := at[t]
		if !ok {
			continue
		}
		if err := r.charge(1, nl, nr); err != nil {
			return nil, err
		}
		out.T = append(out.T, t)
		out.V = append(out.V, f(a.V[i], bv))
	}
	return out, nil
}

// pairPoints is the points of a pair of items, when either is a series.
func (r *Run) pairPoints(a, b Item, f func(x, y float64) float64, nl, nr int) (*Samples, error) {
	switch {
	case a.Pts != nil && b.Pts != nil:
		return r.seriesSeries(a.Pts, b.Pts, f, nl, nr)
	case a.Pts != nil:
		return r.seriesNumber(a.Pts, b.V, false, f, nl, nr)
	default:
		return r.seriesNumber(b.Pts, a.V, true, f, nl, nr)
	}
}
