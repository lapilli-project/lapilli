package replaydiff

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"sort"
	"strconv"
	"time"

	"github.com/prometheus/prometheus/model/histogram"
	"github.com/prometheus/prometheus/model/labels"
	"github.com/prometheus/prometheus/model/value"
	"github.com/prometheus/prometheus/promql"
	"github.com/prometheus/prometheus/promql/parser"
	"github.com/prometheus/prometheus/storage"
	"github.com/prometheus/prometheus/tsdb/chunkenc"
	"github.com/prometheus/prometheus/tsdb/chunks"
	"github.com/prometheus/prometheus/util/annotations"
)

// Series is one made-up series: a value at each sample time, absent where
// Missing says.
type Series struct {
	Labels labels.Labels
	Values []float64
	// Missing are the samples the series doesn't have. The first of a run of
	// them is a staleness marker, as a scrape that no longer finds a series
	// leaves, when the series had a sample before it.
	Missing []bool
}

// Data is the series a rule is given: samples every Every from Start.
type Data struct {
	Start  time.Time
	Every  time.Duration
	Series []Series
}

type sample struct {
	t int64
	f float64
}

func (s sample) T() int64                      { return s.t }
func (s sample) ST() int64                     { return 0 }
func (s sample) F() float64                    { return s.f }
func (s sample) H() *histogram.Histogram       { return nil }
func (s sample) FH() *histogram.FloatHistogram { return nil }
func (s sample) Type() chunkenc.ValueType      { return chunkenc.ValFloat }
func (s sample) Copy() chunks.Sample           { return s }

// stale reports whether sample i of s is where it goes stale.
func (s Series) stale(i int) bool { return s.Missing[i] && i > 0 && !s.Missing[i-1] }

// Querier gives Prometheus's engine the series, as its storage would.
func (d *Data) Querier(mint, maxt int64) (storage.Querier, error) {
	return &querier{d, mint, maxt}, nil
}

type querier struct {
	d          *Data
	mint, maxt int64
}

func (q *querier) Select(_ context.Context, sorted bool, hints *storage.SelectHints, ms ...*labels.Matcher) storage.SeriesSet {
	mint, maxt := q.mint, q.maxt
	if hints != nil && hints.Start != 0 {
		mint, maxt = hints.Start, hints.End
	}
	var out []storage.Series
series:
	for _, s := range q.d.Series {
		for _, m := range ms {
			if !m.Matches(s.Labels.Get(m.Name)) {
				continue series
			}
		}
		every := q.d.Every.Milliseconds()
		start := q.d.Start.UnixMilli()
		i := 0
		if mint > start {
			i = int((mint - start + every - 1) / every)
		}
		var smp []chunks.Sample
		for ; i < len(s.Values) && start+int64(i)*every <= maxt; i++ {
			switch {
			case !s.Missing[i]:
				smp = append(smp, sample{start + int64(i)*every, s.Values[i]})
			case s.stale(i):
				smp = append(smp, sample{start + int64(i)*every, math.Float64frombits(value.StaleNaN)})
			}
		}
		if len(smp) > 0 {
			out = append(out, storage.NewListSeries(s.Labels, smp))
		}
	}
	if sorted {
		sort.Slice(out, func(i, j int) bool { return labels.Compare(out[i].Labels(), out[j].Labels()) < 0 })
	}
	return &seriesSet{series: out}
}

func (q *querier) LabelValues(context.Context, string, *storage.LabelHints, ...*labels.Matcher) ([]string, annotations.Annotations, error) {
	return nil, nil, nil
}

func (q *querier) LabelNames(context.Context, *storage.LabelHints, ...*labels.Matcher) ([]string, annotations.Annotations, error) {
	return nil, nil, nil
}

func (q *querier) Close() error { return nil }

type seriesSet struct {
	series []storage.Series
	at     int
}

func (s *seriesSet) Next() bool                        { s.at++; return s.at <= len(s.series) }
func (s *seriesSet) At() storage.Series                { return s.series[s.at-1] }
func (s *seriesSet) Err() error                        { return nil }
func (s *seriesSet) Warnings() annotations.Annotations { return nil }

var promParser = parser.NewParser(parser.Options{})

// engine is Prometheus's, as a server runs it with its defaults: subqueries
// without a step take the evaluation interval.
func engine(every time.Duration) *promql.Engine {
	return promql.NewEngine(promql.EngineOpts{
		MaxSamples: 50_000_000, Timeout: time.Minute, LookbackDelta: 5 * time.Minute,
		EnableAtModifier: true, EnableNegativeOffset: true, Parser: promParser,
		NoStepSubqueryIntervalFn: func(int64) int64 { return every.Milliseconds() },
	})
}

// Range is Prometheus's answer to a range query over the data.
func (d *Data) Range(ctx context.Context, e *promql.Engine, expr string, start, end time.Time, step time.Duration) (promql.Matrix, error) {
	q, err := e.NewRangeQuery(ctx, d, nil, expr, start, end, step)
	if err != nil {
		return nil, err
	}
	res := q.Exec(ctx)
	if res.Err != nil {
		q.Close()
		return nil, res.Err
	}
	m, err := res.Matrix()
	if err != nil {
		q.Close()
		return nil, err
	}
	out := make(promql.Matrix, len(m))
	for i, s := range m {
		out[i] = promql.Series{Metric: s.Metric.Copy(), Floats: append([]promql.FPoint(nil), s.Floats...)}
	}
	q.Close()
	return out, nil
}

// API serves the data as Prometheus's /api/v1/query_range does, which is
// what Lapilli's replay asks.
func (d *Data) API(every time.Duration) http.Handler {
	e := engine(every)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/query_range" {
			http.NotFound(w, r)
			return
		}
		seconds := func(s string) time.Time {
			f, _ := strconv.ParseFloat(s, 64)
			return time.UnixMilli(int64(math.Round(f * 1000))).UTC()
		}
		step, err := strconv.ParseFloat(r.FormValue("step"), 64)
		if err != nil {
			dur, err := time.ParseDuration(r.FormValue("step"))
			if err != nil {
				http.Error(w, "step", http.StatusBadRequest)
				return
			}
			step = dur.Seconds()
		}
		m, err := d.Range(r.Context(), e, r.FormValue("query"), seconds(r.FormValue("start")), seconds(r.FormValue("end")),
			time.Duration(step*float64(time.Second)))
		w.Header().Set("Content-Type", "application/json")
		if err != nil {
			w.WriteHeader(http.StatusUnprocessableEntity)
			json.NewEncoder(w).Encode(map[string]any{"status": "error", "errorType": "execution", "error": err.Error()})
			return
		}
		type result struct {
			Metric map[string]string `json:"metric"`
			Values [][2]any          `json:"values"`
		}
		out := []result{}
		for _, s := range m {
			res := result{Metric: s.Metric.Map(), Values: make([][2]any, len(s.Floats))}
			for i, p := range s.Floats {
				res.Values[i] = [2]any{float64(p.T) / 1000, strconv.FormatFloat(p.F, 'f', -1, 64)}
			}
			out = append(out, res)
		}
		json.NewEncoder(w).Encode(map[string]any{"status": "success", "data": map[string]any{"resultType": "matrix", "result": out}})
	})
}
