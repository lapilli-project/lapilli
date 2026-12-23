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

// changed is errorsRule with another threshold or "for".
func changed(t *testing.T, query, past, pending string) rules.Rule {
	t.Helper()
	rs, err := rules.Parse([]byte(`apiVersion: 1
groups:
  - name: shop
    folder: Ops
    interval: 1m
    rules:
      - uid: errors
        title: Errors
        condition: C
        for: ` + pending + `
        data:
          - {refId: A, datasourceUid: es, relativeTimeRange: {from: 300, to: 0}, model: {refId: A, query: "` + query + `", metrics: [{id: "1", type: count}], bucketAggs: [{id: "2", type: date_histogram, settings: {interval: 1m}}]}}
          - {refId: B, datasourceUid: __expr__, model: {refId: B, type: reduce, expression: A, reducer: sum}}
          - {refId: C, datasourceUid: __expr__, model: {refId: C, type: threshold, expression: B, conditions: [{evaluator: {type: gt, params: [` + past + `]}}]}}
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

// Two sides of a comparison replayed at once search what they ask alike once,
// and take it from the run's cap once.
func TestSearchSharedBetweenSides(t *testing.T) {
	was := changed(t, "status:500", "5", "0s")
	// sides replays was beside is with a cap of most evaluations, and says
	// what was asked, and each side's firings and reason.
	sides := func(is rules.Rule, most, perRule, parallel int) (int, [2]int, [2]string) {
		t.Helper()
		f := &fakeSearcher{answer: quiet}
		ctx := WithSearches(context.Background(), NewSearches(f, most, perRule, 0))
		ran, fired := RunEach(ctx, nil, [][]Version{{{Rules: []rules.Rule{was}}}, {{Rules: []rules.Rule{is}}}},
			searchFrom, searchFrom.Add(time.Hour), time.Minute, parallel)
		return f.asked, [2]int{len(fired[0]), len(fired[1])}, [2]string{ran[0][0].Unsupported, ran[1][0].Unsupported}
	}
	one, _, _ := sides(was, 10_000, 10_000, 1)
	if one == 0 {
		t.Fatal("nothing asked")
	}
	longer := changed(t, "status:500", "5", "5m")
	f := &fakeSearcher{answer: quiet}
	Run(WithSearches(context.Background(), NewSearches(f, 10_000, 10_000, 0)), nil, []Version{{Rules: []rules.Rule{longer}}},
		searchFrom, searchFrom.Add(time.Hour), time.Minute, 1)
	lookingBack := f.asked
	if lookingBack <= one {
		t.Fatalf("a longer \"for\" asks %d, the rule %d", lookingBack, one)
	}
	for _, c := range []struct {
		name  string
		is    rules.Rule
		asked int
		fires [2]int
	}{
		{"another threshold", changed(t, "status:500", "100", "0s"), one, [2]int{1, 0}},
		{"a longer for", longer, lookingBack, [2]int{1, 1}},
		{"another query", changed(t, "status:503", "5", "0s"), 2 * one, [2]int{1, 1}},
	} {
		for _, parallel := range []int{1, 4} {
			// The cap is exactly what is asked: nothing is counted twice.
			asked, fires, why := sides(c.is, c.asked, 10_000, parallel)
			if asked != c.asked || fires != c.fires || why != [2]string{} {
				t.Errorf("%s, parallel %d: asked %d of %d, fired %v, %q", c.name, parallel, asked, c.asked, fires, why)
			}
		}
	}
	// Each rule's own total is what --grafana-searches-per-rule holds.
	asked, _, why := sides(changed(t, "status:500", "100", "0s"), 10_000, one-1, 1)
	if asked != 0 || !strings.Contains(why[0], "per-rule") || !strings.Contains(why[1], "per-rule") {
		t.Error(asked, why)
	}
}

// stuckSearcher is a Searcher whose first search waits for release, and then fails
// with err.
type stuckSearcher struct {
	fakeSearcher
	once             sync.Once
	entered, release chan struct{}
	err              error
	mu               sync.Mutex
	calls            int
}

func (h *stuckSearcher) Search(ctx context.Context, q rules.Search, windows []SearchWindow, got func(int, SearchAnswer) error) error {
	h.mu.Lock()
	h.calls++
	h.mu.Unlock()
	var err error
	if q.UID == "es" {
		h.once.Do(func() {
			close(h.entered)
			<-h.release
			err = h.err
		})
	}
	if err != nil {
		return err
	}
	return h.fakeSearcher.Search(ctx, q, windows, got)
}

// waiting is a context that says when something waits on it.
type waiting struct {
	context.Context
	once *sync.Once
	on   chan struct{}
}

func (w waiting) Done() <-chan struct{} {
	w.once.Do(func() { close(w.on) })
	return w.Context.Done()
}

func TestSearchWaitsForTheSameQuery(t *testing.T) {
	q := rules.Search{UID: "es", Type: rules.KindElasticsearch, Model: map[string]any{"query": "a"}}
	asks := []rules.Ask{{Fn: "sum", Searched: true}}
	windows := []SearchWindow{{searchFrom, searchFrom.Add(time.Minute)}, {searchFrom.Add(time.Minute), searchFrom.Add(2 * time.Minute)}}
	type result struct {
		got []searched
		err error
	}
	// both starts two askings of q, the second once the first is in
	// flight, and returns once the second waits for it.
	both := func(err error, most int, second context.Context) (*stuckSearcher, *Searches, chan result, chan result) {
		h := &stuckSearcher{entered: make(chan struct{}), release: make(chan struct{}), err: err}
		h.answer = func(time.Time) SearchAnswer { return documents(1) }
		s := NewSearches(h, most, most, 0)
		ask := func(ctx context.Context, out chan result) {
			got, err := s.fetch(ctx, q, asks, windows)
			out <- result{got, err}
		}
		a, b := make(chan result, 1), make(chan result, 1)
		go ask(context.Background(), a)
		<-h.entered
		w := waiting{second, &sync.Once{}, make(chan struct{})}
		go ask(w, b)
		<-w.on
		return h, s, a, b
	}

	h, s, a, b := both(nil, 2, context.Background())
	// Another query isn't held up meanwhile.
	other := q
	other.UID = "other"
	s.left += len(windows)
	if _, err := s.fetch(context.Background(), other, asks, windows); err != nil {
		t.Fatal(err)
	}
	close(h.release)
	first, then := <-a, <-b
	if first.err != nil || then.err != nil || h.calls != 2 || len(then.got) != 2 || !then.got[0].documents || len(then.got[0].sets[0]) != 1 || s.left != 0 {
		t.Error(first.err, then.err, h.calls, then.got, s.left)
	}

	// The first fails: the second asks itself, and doesn't take its error.
	h, _, a, b = both(errors.New("no such field"), 4, context.Background())
	close(h.release)
	first, then = <-a, <-b
	if first.err == nil || then.err != nil || h.calls != 2 || len(then.got) != 2 || !then.got[0].documents {
		t.Error(first.err, then.err, h.calls, then.got)
	}
	// Within the cap: with none left, it is left out too.
	h, _, a, b = both(errors.New("no such field"), 2, context.Background())
	close(h.release)
	first, then = <-a, <-b
	if first.err == nil || then.err == nil || !strings.Contains(then.err.Error(), "was spent") || h.calls != 1 {
		t.Error(first.err, then.err, h.calls)
	}

	// Cancelled while waiting: it goes, and the first goes on.
	ctx, cancel := context.WithCancel(context.Background())
	h, _, a, b = both(nil, 2, ctx)
	cancel()
	if then = <-b; !errors.Is(then.err, context.Canceled) {
		t.Error(then.err)
	}
	close(h.release)
	if first = <-a; first.err != nil || h.calls != 1 {
		t.Error(first.err, h.calls)
	}
}
