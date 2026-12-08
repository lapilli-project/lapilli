package replay

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"lapilli.dev/internal/prom"
	"lapilli.dev/internal/rules"
)

// lokiStepRule is lokiReduceRule with the query's step set in its model,
// not left to Grafana's intervalMs.
func lokiStepRule(t *testing.T, window int, extra string) rules.Rule {
	t.Helper()
	doc := strings.Replace(lokiReduceDoc(window, extra, "max", 6), "intervalMs: 1000, ", "", 1)
	rs, err := rules.Parse([]byte(doc))
	if err != nil {
		t.Fatal(err)
	}
	rules.Replaying{Kinds: map[string]string{"lk": rules.KindLoki}}.Apply(rs)
	if rs[0].Unsupported != "" || rs[0].Logs != "lk" {
		t.Fatalf("%q %q", rs[0].Unsupported, rs[0].Logs)
	}
	return rs[0]
}

// A Grafana rule that reduces a LogQL query's points under a minute's step
// is asked a batch at a time, each batch with its window in one request
// where a request holds them, and Plan counts what Run sends, by window,
// step, evaluation step and where the group sits in its interval.
func TestPlanLogReduceUnderAMinute(t *testing.T) {
	to := time.Date(2026, 11, 16, 12, 0, 0, 0, time.UTC)
	from := to.Add(-2 * 24 * time.Hour)
	for _, extra := range []string{"", ", step: 15s", ", step: 7s", ", step: 1m"} {
		for _, window := range []int{60, 300, 600, 7200, 10800} {
			for _, step := range []time.Duration{time.Minute, 30 * time.Second} {
				for _, phase := range []time.Duration{0, 17 * time.Second} {
					r := lokiStepRule(t, window, extra)
					r.Phase = phase
					mu := &sync.Mutex{}
					loki := &tallied{mu: mu, name: "grafana/" + r.Logs, by: map[string]int{}, asks: map[request]int{}, loki: true}
					h := WithLogs(noPrometheus{}, func(rules.Rule) (History, error) { return loki, nil })
					vs := []Version{{Rules: []rules.Rule{r}}}
					plan := Plan(h, vs, from, to, step)
					Run(context.Background(), h, vs, from, to, step, 1)
					sent := loki.by[loki.name]
					name := fmt.Sprintf("%q window %ds step %s phase %s", extra, window, step, phase)
					if sent == 0 || plan.Requests != sent || plan.By[loki.name] != sent {
						t.Errorf("%s: Plan counts %d (%v), Run sent %d", name, plan.Requests, plan.By, sent)
					}
					// Where the window and a batch's evaluations fit in a
					// request, each range is one.
					res := time.Second
					if extra != "" {
						res = map[string]time.Duration{", step: 15s": 15 * time.Second, ", step: 7s": 7 * time.Second, ", step: 1m": time.Minute}[extra]
					}
					if res >= time.Minute || int64(time.Duration(window)*time.Second/res)+2 >= prom.LokiRequestSteps(res) {
						continue
					}
					for req := range loki.asks {
						if n := len(prom.Pieces(time.UnixMilli(req.start), time.UnixMilli(req.end), time.Duration(req.step), true)); n != 1 {
							t.Errorf("%s: a range of [%d, %d] is %d requests, want 1", name, req.start, req.end, n)
						}
					}
				}
			}
		}
	}
}

// The requests of a one-second reduce, about 70 a day of replay when a
// batch was cut into pieces of 1,440 points, are one a batch now.
func TestLogReduceRequestsAtASecond(t *testing.T) {
	to := time.Date(2026, 11, 16, 0, 0, 0, 0, time.UTC)
	from := to.Add(-7 * 24 * time.Hour)
	for _, window := range []int{300, 600} {
		r := lokiReduceRule(t, window, "", "max", 10)
		now := Plan(logsOf(&tallied{mu: &sync.Mutex{}, name: "grafana/lk", by: map[string]int{}, asks: map[request]int{}, loki: true}),
			[]Version{{Rules: []rules.Rule{r}}}, from, to, time.Minute).Requests
		// What Run sent before: each batch of 10,000 points cut at 1,440.
		batchesByWindow = false
		var then int
		h := logsOf(cut{pieceCount{&then}, piecesBefore})
		Run(context.Background(), h, []Version{{Rules: []rules.Rule{r}}}, from, to, time.Minute, 1)
		batchesByWindow = true
		t.Logf("window %ds: %d requests in 7 days before, %d now", window, then, now)
		if now*5 > then {
			t.Errorf("window %ds: %d requests, from %d: want under a fifth", window, now, then)
		}
	}
}

// pieceCount answers every range with a point at each step, and counts it.
type pieceCount struct{ n *int }

func (p pieceCount) QueryRange(_ context.Context, _ string, start, end time.Time, step time.Duration) ([]prom.Series, error) {
	*p.n++
	s := prom.Series{Labels: map[string]string{"job": "a"}}
	for t := start; !t.After(end); t = t.Add(step) {
		s.Samples = append(s.Samples, prom.Sample{T: t, V: 1})
	}
	return []prom.Series{s}, nil
}

// sinePoints is a Loki's points for a stand-in: a value at each step from the
// start, from the time alone, with gaps, so that any way of cutting a range
// into requests gives the same points.
type sinePoints struct{ n *atomic.Int64 }

func waveAt(t time.Time) (float64, bool) {
	s := t.Unix()
	return float64((s / 7) % 13), s%97 >= 3
}

func (w sinePoints) QueryRange(_ context.Context, _ string, start, end time.Time, step time.Duration) ([]prom.Series, error) {
	if w.n != nil {
		w.n.Add(1)
	}
	s := prom.Series{Labels: map[string]string{"app": "shop"}}
	for t := start; !t.After(end); t = t.Add(step) {
		if v, ok := waveAt(t); ok {
			s.Samples = append(s.Samples, prom.Sample{T: t, V: v})
		}
	}
	return []prom.Series{s}, nil
}

// cut is a client that sends a range in the pieces by gives, as the Loki
// client does, and joins the answers.
type cut struct {
	h  History
	by func(start, end time.Time, step time.Duration) [][2]time.Time
}

func (c cut) QueryRange(ctx context.Context, expr string, start, end time.Time, step time.Duration) ([]prom.Series, error) {
	var out []prom.Series
	for _, p := range c.by(start, end, step) {
		part, err := c.h.QueryRange(ctx, expr, p[0], p[1], step)
		if err != nil {
			return nil, err
		}
		for _, s := range part {
			found := false
			for i := range out {
				if reflect.DeepEqual(out[i].Labels, s.Labels) {
					out[i].Samples = append(out[i].Samples, s.Samples...)
					found = true
				}
			}
			if !found {
				out = append(out, s)
			}
		}
	}
	return out, nil
}

// piecesBefore are the pieces a Loki's range was cut into when a request
// held 1,440 steps, or as many as its 11,000 points at a finer step.
func piecesBefore(start, end time.Time, step time.Duration) [][2]time.Time {
	chunk := step * 1440
	ms, off := step.Milliseconds(), ((start.UnixMilli()%step.Milliseconds())+step.Milliseconds())%step.Milliseconds()
	g := ms
	for off != 0 {
		g, off = off, g%off
	}
	if n := int64(10000 * g / ms); n >= 1 && n < 1440 {
		chunk = step * time.Duration(n)
	}
	var out [][2]time.Time
	for from := start; !from.After(end); from = from.Add(chunk + step) {
		to := from.Add(chunk)
		if to.After(end) {
			to = end
		}
		out = append(out, [2]time.Time{from, to})
	}
	return out
}

func logsOf(h History) History {
	return WithLogs(noPrometheus{}, func(rules.Rule) (History, error) { return h, nil })
}

// The replay is what it was: every evaluation's result of a rule reading
// LogQL under a minute's step, asked in requests of 10,000 points, is the
// result of asking in requests of 1,440, over a period crossing midnight
// UTC and with a group placed off its step's grid.
func TestLogRequestSizeKeepsTheReplay(t *testing.T) {
	ctx := context.Background()
	day := time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC)
	type try struct {
		name     string
		rule     rules.Rule
		from, to time.Time
		step     time.Duration
	}
	var tries []try
	for _, phase := range []time.Duration{0, 17 * time.Second} {
		for _, window := range []int{300, 600} {
			r := lokiReduceRule(t, window, "", "max", 6)
			r.Phase = phase
			tries = append(tries, try{fmt.Sprintf("grafana 1s window %ds phase %s", window, phase), r, day.Add(-90 * time.Minute), day.Add(150 * time.Minute), time.Minute})
		}
	}
	r15 := lokiStepRule(t, 600, ", step: 15s")
	r15.Phase = 17 * time.Second
	tries = append(tries, try{"grafana 15s phase 17s", r15, day.Add(-6 * time.Hour), day.Add(6 * time.Hour), time.Minute})
	// A Loki ruler's rule evaluated every 30s, placed off the grid of its
	// step: a chunk of the replay is 1,440 of its steps, so its requests
	// are as many before as now.
	ruler := rules.Rule{Name: "R", Group: "g", Logs: rules.LokiRuler, Expr: `sum(rate({app="shop"}[1m])) > 5`, Interval: 30 * time.Second, Phase: 7 * time.Second}
	tries = append(tries, try{"ruler 30s phase 7s", ruler, day.Add(-20 * time.Hour), day.Add(18 * time.Hour), 30 * time.Second})
	for _, c := range tries {
		run := func(by func(start, end time.Time, step time.Duration) [][2]time.Time, before bool) (map[string]any, int64) {
			batchesByWindow = !before
			defer func() { batchesByWindow = true }()
			var n atomic.Int64
			h := logsOf(cut{sinePoints{&n}, by})
			vs := []Version{{Rules: []rules.Rule{c.rule}}}
			series, err := condition(ctx, h, c.rule, c.from, c.to, c.step, true, false)
			if err != nil {
				t.Fatal(c.name, err)
			}
			_, fs := Run(ctx, h, vs, c.from, c.to, c.step, 1)
			return map[string]any{"values": series, "firings": spans(fs)}, n.Load()
		}
		old, nOld := run(piecesBefore, true)
		now, nNow := run(func(s, e time.Time, st time.Duration) [][2]time.Time { return prom.Pieces(s, e, st, true) }, false)
		held := 0
		for _, s := range now["values"].([]prom.Series) {
			held += len(s.Samples)
		}
		if held == 0 {
			t.Errorf("%s: the condition held nowhere: nothing is compared", c.name)
		}
		if !reflect.DeepEqual(old, now) {
			t.Errorf("%s: the replay differs between requests of 1,440 points and of 10,000:\n before %v\n now    %v", c.name, old["firings"], now["firings"])
		}
		t.Logf("%s: %d requests before, %d now, %d evaluations held", c.name, nOld, nNow, held)
		if nNow > nOld || (c.rule.Graph != nil && nNow >= nOld) {
			t.Errorf("%s: %d requests now, from %d", c.name, nNow, nOld)
		}
	}
}

// bigLoki is a Loki that refuses a request of more than limit points as too
// large (its series limit, as it words it), and answers the others with the
// points of sinePoints, on its grid of multiples of the step.
type bigLoki struct {
	limit           int
	served, refused atomic.Int64
	mostServed      atomic.Int64
}

func (l *bigLoki) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	start, _ := strconv.ParseFloat(q.Get("start"), 64)
	end, _ := strconv.ParseFloat(q.Get("end"), 64)
	step, _ := strconv.ParseFloat(q.Get("step"), 64)
	if n := int((end-start)/step) + 1; n > l.limit {
		l.refused.Add(1)
		w.WriteHeader(http.StatusBadRequest)
		fmt.Fprint(w, "maximum number of series (500) reached for a single query; consider reducing the time range")
		return
	} else if int64(n) > l.mostServed.Load() {
		l.mostServed.Store(int64(n))
	}
	l.served.Add(1)
	ms := int64(step * 1000)
	var vals []string
	for p := (int64(start*1000) / ms) * ms; p <= int64(end*1000); p += ms {
		if v, ok := waveAt(time.UnixMilli(p)); ok {
			vals = append(vals, fmt.Sprintf(`[%s,"%g"]`, strconv.FormatFloat(float64(p)/1000, 'f', -1, 64), v))
		}
	}
	fmt.Fprintf(w, `{"status":"success","data":{"resultType":"matrix","result":[{"metric":{"app":"shop"},"values":[%s]}]}}`, strings.Join(vals, ","))
}

// A request of 10,000 points whose answer a Loki refuses as too large is
// halved until it is taken, and the replay is what it is when the requests
// are of 1,440 points: a rule that could be backtested still can.
func TestLogRequestTooLargeIsHalved(t *testing.T) {
	ctx := context.Background()
	day := time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC)
	from, to := day.Add(-time.Hour), day.Add(time.Hour)
	r := lokiReduceRule(t, 600, "", "max", 6)
	replay := func(limit int, before bool) ([]prom.Series, *bigLoki) {
		batchesByWindow = !before
		defer func() { batchesByWindow = true }()
		l := &bigLoki{limit: limit}
		srv := httptest.NewServer(l)
		defer srv.Close()
		h := logsOf(prom.New(srv.URL, "test", prom.Loki()))
		if before {
			h = logsOf(cut{prom.New(srv.URL, "test", prom.Loki()), piecesBefore})
		}
		series, err := condition(ctx, h, r, from, to, time.Minute, true, false)
		if err != nil {
			t.Fatal(err)
		}
		return series, l
	}
	// Loki takes 1,500 points: every request of the old size is taken.
	want, small := replay(1500, true)
	if small.refused.Load() != 0 || len(want) == 0 {
		t.Fatalf("the old size: %d refused, %d series", small.refused.Load(), len(want))
	}
	got, big := replay(1500, false)
	if big.refused.Load() == 0 {
		t.Fatal("no request was refused as too large: the halving is not tried")
	}
	if big.mostServed.Load() > 1500 {
		t.Errorf("a request of %d points was served over the limit of 1,500", big.mostServed.Load())
	}
	if !reflect.DeepEqual(want, got) {
		t.Errorf("the replay differs when requests of 10,000 points are halved to what Loki takes")
	}
	t.Logf("%d requests served and %d refused, against %d requests of the old size", big.served.Load(), big.refused.Load(), small.served.Load())
}
