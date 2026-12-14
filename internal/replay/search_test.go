package replay

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"lapilli.dev/internal/rules"
)

// fakeSearcher answers each window as answer says, counting the evaluations
// asked.
type fakeSearcher struct {
	mu     sync.Mutex
	asked  int
	answer func(end time.Time) SearchAnswer
	err    error
}

func (f *fakeSearcher) Search(_ context.Context, _ rules.Search, windows []SearchWindow, got func(int, SearchAnswer) error) error {
	if f.err != nil {
		return f.err
	}
	for i, w := range windows {
		f.mu.Lock()
		f.asked++
		f.mu.Unlock()
		if err := got(i, f.answer(w.To)); err != nil {
			return err
		}
	}
	return nil
}

var searchFrom = time.Date(2026, 11, 2, 0, 0, 0, 0, time.UTC)

// errorsRule is a rule of a count over five minutes, summed, past 5.
func errorsRule(t *testing.T, title, query string) rules.Rule {
	t.Helper()
	rs, err := rules.Parse([]byte(`apiVersion: 1
groups:
  - name: shop
    folder: Ops
    interval: 1m
    rules:
      - uid: ` + strings.ToLower(title) + `
        title: ` + title + `
        condition: C
        for: 0s
        data:
          - {refId: A, datasourceUid: es, relativeTimeRange: {from: 300, to: 0}, model: {refId: A, query: "` + query + `", metrics: [{id: "1", type: count}], bucketAggs: [{id: "2", type: date_histogram, settings: {interval: 1m}}]}}
          - {refId: B, datasourceUid: __expr__, model: {refId: B, type: reduce, expression: A, reducer: sum}}
          - {refId: C, datasourceUid: __expr__, model: {refId: C, type: threshold, expression: B, conditions: [{evaluator: {type: gt, params: [5]}}]}}
`))
	if err != nil {
		t.Fatal(err)
	}
	rules.Replaying{Searches: true, Kinds: map[string]string{"es": rules.KindElasticsearch}}.Apply(rs)
	if rs[0].Unsupported != "" {
		t.Fatal(rs[0].Unsupported)
	}
	return rs[0]
}

func documents(v float64) SearchAnswer {
	return SearchAnswer{Series: []SearchSeries{{Labels: map[string]string{}, Values: []float64{v}}}, Documents: true}
}

// quiet has documents all along, 10 of them in the windows ending from the
// 30th to the 39th minute.
func quiet(end time.Time) SearchAnswer {
	if d := end.Sub(searchFrom); d >= 30*time.Minute && d < 40*time.Minute {
		return documents(10)
	}
	return documents(1)
}

func TestSearchReplay(t *testing.T) {
	r := errorsRule(t, "Errors", "status:500")
	f := &fakeSearcher{answer: quiet}
	ctx := WithSearches(context.Background(), NewSearches(f, 1000, 1000, 0))
	replayed := func(ctx context.Context, rs ...rules.Rule) ([]rules.Rule, int, []string) {
		known, fs := Run(ctx, nil, []Version{{Rules: rs}}, searchFrom, searchFrom.Add(time.Hour), time.Minute, 2)
		var said []string
		for _, x := range fs {
			said = append(said, x.Rule+" "+x.Start.Sub(searchFrom).String()+" "+x.End.Sub(searchFrom).String())
		}
		return known, len(fs), said
	}
	known, n, said := replayed(ctx, r)
	if known[0].Unsupported != "" || n != 1 || !strings.HasPrefix(said[0], "Errors 30m0s ") {
		t.Fatal(known[0].Unsupported, said)
	}
	// Asked again, as a near miss asks, it is read back.
	asked := f.asked
	if asked == 0 {
		t.Fatal("nothing asked")
	}
	if _, n2, _ := replayed(ctx, r); n2 != 1 || f.asked != asked {
		t.Errorf("asked %d, then %d", asked, f.asked)
	}

	// A rule past the cap of one rule is left out whole, and asks nothing.
	f = &fakeSearcher{answer: quiet}
	known, n, _ = replayed(WithSearches(context.Background(), NewSearches(f, 1000, 10, 0)), r)
	if n != 0 || f.asked != 0 || !strings.HasPrefix(known[0].Unsupported, rules.SearchLeftOut) || !strings.Contains(known[0].Unsupported, "past --grafana-searches-per-rule 10") {
		t.Error(n, f.asked, known[0].Unsupported)
	}
	if !known[0].FromHistory() {
		t.Error("a rule left out is judged from Grafana's history")
	}

	// The run's cap goes to the rules that ask least first, then by name.
	f = &fakeSearcher{answer: quiet}
	known, _, _ = replayed(WithSearches(context.Background(), NewSearches(f, 70, 1000, 0)), errorsRule(t, "Zz", "a"), errorsRule(t, "Aa", "b"))
	left := map[string]string{}
	for _, k := range known {
		left[k.Name] = k.Unsupported
	}
	if left["Aa"] != "" || !strings.Contains(left["Zz"], "the run's --grafana-searches 70 was spent") {
		t.Errorf("%q", left)
	}

	// No searcher, or a search that fails: left out, with why.
	known, n, _ = replayed(context.Background(), r)
	if n != 0 || !strings.Contains(known[0].Unsupported, "there is no Grafana to search") {
		t.Error(n, known[0].Unsupported)
	}
	f = &fakeSearcher{err: errors.New("the search failed (HTTP 400): no such field")}
	known, n, _ = replayed(WithSearches(context.Background(), NewSearches(f, 1000, 1000, 0)), r)
	if n != 0 || !strings.HasPrefix(known[0].Unsupported, rules.SearchLeftOut) || !strings.Contains(known[0].Unsupported, "no such field") {
		t.Error(n, known[0].Unsupported)
	}
}

// An empty window is NoData only of a query seen to hold documents: before
// then, no data and no history can't be told apart.
func TestSearchNoData(t *testing.T) {
	r := errorsRule(t, "Errors", "status:500")
	run := func(answer func(time.Time) SearchAnswer) []string {
		ctx := WithSearches(context.Background(), NewSearches(&fakeSearcher{answer: answer}, 10_000, 10_000, 0))
		known, fs := Run(ctx, nil, []Version{{Rules: []rules.Rule{r}}}, searchFrom, searchFrom.Add(time.Hour), time.Minute, 1)
		if known[0].Unsupported != "" {
			t.Fatal(known[0].Unsupported)
		}
		var said []string
		for _, x := range fs {
			said = append(said, x.Rule+" "+x.Start.Sub(searchFrom).String())
		}
		return said
	}
	if got := run(func(time.Time) SearchAnswer { return SearchAnswer{} }); len(got) != 0 {
		t.Errorf("an index never seen to hold anything: %v", got)
	}
	// Documents the day before, then none.
	got := run(func(end time.Time) SearchAnswer {
		if end.Before(searchFrom) {
			return documents(1)
		}
		return SearchAnswer{}
	})
	if len(got) != 1 {
		t.Errorf("seen, then nothing: %v", got)
	}
}

// What is counted without asking is what a replay asks.
func TestSearchPlan(t *testing.T) {
	r := errorsRule(t, "Errors", "status:500")
	to := searchFrom.Add(time.Hour)
	f := &fakeSearcher{answer: quiet}
	Run(WithSearches(context.Background(), NewSearches(f, 1000, 1000, 0)), nil, []Version{{Rules: []rules.Rule{r}}}, searchFrom, to, time.Minute, 1)
	if p := Plan(nil, []Version{{Rules: []rules.Rule{r}}}, searchFrom, to, time.Minute); p.By["grafana/es"] != f.asked || p.Requests != f.asked {
		t.Errorf("planned %v, asked %d", p.By, f.asked)
	}
	plans := SearchPlans([]rules.Rule{r}, searchFrom, to, time.Minute, 1000, 1000)
	if len(plans) != 1 || plans[0].Evaluations != f.asked || plans[0].LeftOut != "" {
		t.Errorf("%+v, asked %d", plans, f.asked)
	}
	if plans = SearchPlans([]rules.Rule{r}, searchFrom, to, time.Minute, 10, 1000); !strings.Contains(plans[0].LeftOut, "--grafana-searches 10 was spent") {
		t.Errorf("%+v", plans)
	}
}

// A copy of a rule with another for reads the run's cache; the numbers
// kept count against --max-samples.
func TestSearchCache(t *testing.T) {
	r := errorsRule(t, "Errors", "status:500")
	f := &fakeSearcher{answer: quiet}
	ctx := WithSearches(context.Background(), NewSearches(f, 1000, 1000, 0))
	run := func(ctx context.Context, r rules.Rule) []rules.Rule {
		known, _ := Run(ctx, nil, []Version{{Rules: []rules.Rule{r}}}, searchFrom, searchFrom.Add(time.Hour), time.Minute, 1)
		return known
	}
	longer := r
	longer.For = 5 * time.Minute
	run(ctx, longer)
	asked := f.asked
	// A shorter for asks nothing more: its evaluations are among those.
	if k := run(ctx, r); k[0].Unsupported != "" || f.asked != asked {
		t.Errorf("%q: asked %d, then %d", k[0].Unsupported, asked, f.asked)
	}
	k := run(WithSearches(context.Background(), NewSearches(&fakeSearcher{answer: quiet}, 1000, 1000, 10)), r)
	if !strings.HasPrefix(k[0].Unsupported, rules.SearchLeftOut) || !strings.Contains(k[0].Unsupported, "--max-samples 10") {
		t.Errorf("%q", k[0].Unsupported)
	}
}

// The probe of the day before asks no more than the rule's cap has left, and
// what a searcher asks again is taken from the run's cap.
func TestSearchCapsBeyondTheEvaluations(t *testing.T) {
	rs, err := rules.Parse([]byte(`apiVersion: 1
groups:
  - name: shop
    folder: Ops
    interval: 1m
    rules:
      - uid: quiet
        title: Quiet
        condition: C
        for: 0s
        data:
          - {refId: A, datasourceUid: es, relativeTimeRange: {from: 10, to: 0}, model: {refId: A, metrics: [{id: "1", type: count}], bucketAggs: [{id: "2", type: date_histogram, settings: {interval: 1s}}]}}
          - {refId: B, datasourceUid: __expr__, model: {refId: B, type: reduce, expression: A, reducer: sum}}
          - {refId: C, datasourceUid: __expr__, model: {refId: C, type: threshold, expression: B, conditions: [{evaluator: {type: lt, params: [1]}}]}}
`))
	if err != nil {
		t.Fatal(err)
	}
	rules.Replaying{Searches: true, Kinds: map[string]string{"es": rules.KindElasticsearch}}.Apply(rs)
	to := searchFrom.Add(time.Hour)
	evaluations := SearchPlans(rs, searchFrom, to, time.Minute, 1_000_000, 1_000_000)[0].Evaluations
	f := &fakeSearcher{answer: func(time.Time) SearchAnswer {
		return SearchAnswer{Series: []SearchSeries{{Values: []float64{0}}}}
	}}
	ctx := WithSearches(context.Background(), NewSearches(f, 1_000_000, evaluations+100, 0))
	k, _ := Run(ctx, nil, []Version{{Rules: rs}}, searchFrom, to, time.Minute, 1)
	if k[0].Unsupported != "" || !k[0].SearchedBare || f.asked > evaluations+100 {
		t.Errorf("%q bare %v: asked %d of %d and 100 more", k[0].Unsupported, k[0].SearchedBare, f.asked, evaluations)
	}

	s := NewSearches(f, 5, 5, 0)
	ctx = WithSearches(context.Background(), s)
	if !ChargeAgain(ctx, 3) || ChargeAgain(ctx, 3) || !ChargeAgain(ctx, 2) || ChargeAgain(ctx, 1) || !ChargeAgain(context.Background(), 1) {
		t.Error("the run's cap holds what is asked again")
	}
}

// A search of no window is left out, not divided by (rules refuses it
// before).
func TestSearchProbeNoWindow(t *testing.T) {
	q := errorsRule(t, "Errors", "status:500").Graph.Searched["A"]
	q.From = q.To
	f := &fakeSearcher{answer: quiet}
	_, err := NewSearches(f, 1000, 1000, 0).searchProbe(context.Background(), q, 0, searchFrom)
	var left *searchLeft
	if !errors.As(err, &left) || f.asked != 0 {
		t.Errorf("%v, %d asked", err, f.asked)
	}
}
